local function f()
    local sum=0
    for i=1,10 do
        local rec={}
        rec.x=i
        rec.y=10
        rec.meta={weight=2}
        sum=sum+rec.x+rec.y+rec.meta.weight
        sum=sum+rec.x+rec.y+rec.meta.weight
    end
    return sum
end
return f()
